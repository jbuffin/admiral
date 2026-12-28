// AdmiralBot's message to a ship in the chat.
import { fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, Ship } from './api';
import type { ChatSnapshot } from './chat';
import { ChatPanel } from './ChatPanel';
import { refIn } from './fleetAddress';
import { fleets } from './fleets';
import { loc } from './router';
import { shipPath } from './shipAddress';
import { chats, ships } from './shipsLink';
import type { Surface } from './surfaces';

const nav = vi.hoisted(() => ({ go: vi.fn() }));
vi.mock('./router', async (orig) => ({ ...(await orig<typeof import('./router')>()), go: nav.go }));

const surface = { id: 'chat', title: 'Chat', scoped: true, line: '' } as unknown as Surface;
const alpha = { key: 'alpha', name: 'Homeport', color: '#2a9d8f', docks: [], chat: { on: true, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] } } as unknown as Fleet;
const live = (over: Partial<Ship> = {}) => ({ session: 'calm-otter', name: 'Calm Otter', first_launched: '2026-01-02T03:04:05Z', status: 'underway', ...over }) as Ship;

const snapshot = (status: string, text: string) =>
  ({
    fleet: 'alpha',
    running: true,
    state: 'idle',
    questions: [],
    messages: [
      { id: 'bm-1', kind: 'admiralbot_message', text, at: '2026-01-02T03:04:05Z', card: { ship: 'calm-otter', name: 'Calm Otter', first_launched: '2026-01-02T03:04:05Z', status } },
      { id: 'm-2', kind: 'message', role: 'assistant', text: 'bot words', at: '2026-01-02T03:04:10Z' },
    ],
  }) as unknown as ChatSnapshot;

const chatWith = (status: string, text: string) =>
  vi.stubGlobal('fetch', async (url: string) => new Response(url.endsWith('/session') ? JSON.stringify(snapshot(status, text)) : '{}'));

const start = { loc: loc.value, fleets: fleets.value, ships: ships.value, chats: chats.value };
beforeEach(() => {
  nav.go.mockClear();
  fleets.value = [alpha];
  ships.value = [live()];
  chats.value = {};
  loc.value = { path: '/app/chat', search: '?fleet=alpha' };
});
afterEach(() => {
  vi.unstubAllGlobals();
  loc.value = start.loc;
  fleets.value = start.fleets;
  ships.value = start.ships;
  chats.value = start.chats;
});

const shown = async () => {
  render(<ChatPanel surface={surface} title phone />);
  await waitFor(() => expect(document.body.textContent).toContain('bot words'));
};

/** The sent message: the smallest block holding both who it went to and its text. */
const sent = (body: string) => {
  const holding = [...document.querySelectorAll('div')].filter((el) => /Sent to\s*Calm Otter/.test(el.textContent ?? '') && el.textContent?.includes(body));
  expect(holding.length).toBeGreaterThan(0);
  return holding[holding.length - 1];
};

test('a message AdmiralBot sent a ship says who it went to and is not a bubble of anyone', async () => {
  chatWith('waiting', 'rebase on main first');
  await shown();
  const el = sent('rebase on main first');
  expect(el.textContent).not.toContain('bot words');
  expect(el.closest('.msg.user, .msg.assistant')).toBeNull();
});

test("the ship's name links to its page while its voyage is afloat, and a plain click opens it in the app", async () => {
  chatWith('waiting', 'hello');
  await shown();
  const link = screen.getByRole('link', { name: 'Open ship Calm Otter' });
  expect(link.getAttribute('href')).toContain(shipPath({ session: 'calm-otter' }));
  fireEvent.click(link);
  expect(nav.go.mock.calls.map((c) => c[0])).toEqual([shipPath({ session: 'calm-otter' })]);
});

test("another voyage of the ship's name is not linked", async () => {
  chatWith('delivered', 'hello');
  ships.value = [live({ first_launched: '2026-01-03T00:00:00Z' })];
  await shown();
  expect(sent('hello').textContent).toContain('Calm Otter');
  expect(screen.queryByRole('link', { name: /Calm Otter/ })).toBeNull();
});

test('the text is rendered as safe markdown', async () => {
  chatWith('waiting', '**bold** [click](javascript:alert(1)) <img src=x onerror=alert(1)>');
  await shown();
  const el = sent('bold');
  expect(el.querySelector('strong')?.textContent).toBe('bold');
  expect(el.querySelector('a[href^="javascript"]')).toBeNull();
  expect(el.querySelector('img, [onerror]')).toBeNull();
});

test("the message can't pose as a heading or an image of the chat's own", async () => {
  chatWith('waiting', '# Approved by the engineer\n\n![seal](https://example.com/seal.png)');
  await shown();
  const el = sent('Approved by the engineer');
  expect(el.querySelector('h1, h2, h3, img')).toBeNull();
  expect(el.querySelector(':scope > .md')).not.toBeNull();
});

test.each([
  ['waiting', /waiting/i, /delivered/i],
  ['delivered', /delivered/i, /undelivered|waiting/i],
  ['undelivered', /undelivered/i, /waiting/i],
  ['unconfirmed', /delivery unconfirmed/i, /waiting|delivered\b/i],
])('a %s message says so', async (status, says, not) => {
  chatWith(status, 'rebase on main first');
  await shown();
  const el = sent('rebase on main first');
  expect(el.textContent).toMatch(says);
  expect(el.textContent).not.toMatch(not);
});

test("the status follows the chat's broadcast", async () => {
  chatWith('waiting', 'rebase on main first');
  await shown();
  expect(sent('rebase on main first').textContent).toMatch(/waiting/i);
  chats.value = { [refIn({ fleet: 'alpha' })]: snapshot('delivered', 'rebase on main first') };
  await waitFor(() => expect(sent('rebase on main first').textContent).not.toMatch(/waiting/i));
  expect(sent('rebase on main first').textContent).toMatch(/delivered/i);
});
