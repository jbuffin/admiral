/** The bridge's Inbox rail: which ship's items it lists, when it shows, and answering in it. */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import * as api from './api';
import type { Ship } from './api';
import { watchAttention } from './attention';
import { HOLD_MS, type InboxItem } from './inbox';
import { STACKED_QUERY } from './InboxPanel';
import { itemApi } from './shipAddress';
import { ShipInboxCue, ShipInboxRail } from './ShipInboxRail';
import { inboxItems, inboxLoaded, ships, shipsLoaded, watchShips } from './shipsLink';

vi.mock('./api', async (orig) => {
  const actual = await orig<typeof import('./api')>();
  return { ...actual, call: vi.fn(actual.call) };
});
const start = { items: inboxItems.value, ships: ships.value, shipsLoaded: shipsLoaded.value, inbox: inboxLoaded.value };

const media = { stacked: false, listeners: new Set<() => void>() };

beforeEach(() => {
  localStorage.clear();
  media.stacked = false;
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')));
  vi.stubGlobal('matchMedia', (query: string) => ({
    get matches() {
      return query === STACKED_QUERY && media.stacked;
    },
    addEventListener: (_: string, fn: () => void) => media.listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => media.listeners.delete(fn),
  }));
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.mocked(api.call).mockClear();
  media.listeners.clear();
  inboxItems.value = start.items;
  ships.value = start.ships;
  shipsLoaded.value = start.shipsLoaded;
  inboxLoaded.value = start.inbox;
});

// The shared inbox queue outlives a test, so each test names its own ships and items.
const shipOf = (session: string, name: string) => ({ session, name, harness: 'codex', status: 'underway', fleet: 'alpha', fleet_color: '#2a9d8f', launched: '2026-01-01T08:00:00Z', crew: [], prs: [] }) as unknown as Ship;

const item = (session: string, id: string, kind: 'question' | 'review', title: string, hour: number) =>
  ({
    id,
    session,
    name: session,
    kind,
    title,
    version: 1,
    created: `2026-01-01T${String(hour).padStart(2, '0')}:00:00Z`,
    ...(kind === 'question' ? { question: { questions: [{ id: 'p', text: title, options: [{ label: '80' }, { label: '8080' }] }] } } : { review: { summary: title } }),
  }) as unknown as InboxItem;

function board(ship: Ship, ...items: InboxItem[]) {
  ships.value = [ship];
  inboxItems.value = items;
  shipsLoaded.value = true;
  inboxLoaded.value = true;
  return render(
    <>
      <ShipInboxRail ship={ship} phone={false} />
      <ShipInboxCue ship={ship} phone={false} />
    </>,
  );
}

// An open ships socket that keeps what the page sends on it.
function shipsSocket() {
  const sent: { type: string }[] = [];
  vi.stubGlobal(
    'WebSocket',
    class {
      readyState = 1;
      send = (m: string) => sent.push(JSON.parse(m));
      close() {}
    },
  );
  return { sent, stop: watchShips() };
}

const rail = () => screen.queryByRole('complementary', { name: 'Inbox' });
const findRail = () => screen.findByRole('complementary', { name: 'Inbox' });
const waitingRow = () => screen.queryByRole('link', { name: /Go to Inbox/ });

test("boarding a ship with an open question shows a rail of that ship's items alone, questions first and then reviews, both newest first", async () => {
  board(
    shipOf('a-own', 'Calm Otter'),
    item('a-own', 'a-q', 'question', 'Which port?', 11),
    item('a-own', 'a-r', 'review', 'Review the diff', 10),
    item('a-other', 'a-b', 'question', 'Another ship asks', 8),
    item('_chat-alpha', 'a-c', 'question', 'AdmiralBot asks', 9),
  );
  const side = await findRail();
  expect(within(side).getByRole('heading', { name: /^Inbox · Calm Otter/ }).textContent).toMatch(/needs an answer newest first.*to review newest first/i);
  const rows = within(side).getAllByRole('listitem');
  expect(rows).toHaveLength(2);
  expect(rows[0].textContent).toContain('Which port?');
  expect(rows[1].textContent).toContain('Review the diff');
  expect(waitingRow()).toBeNull();
});

test('a question is answered in the rail through its Inbox answer route, folds there, and the rail leaves after the hold', async () => {
  const socket = shipsSocket();
  try {
    board(shipOf('b-own', 'Brisk Heron'), item('b-own', 'b-r', 'review', 'Review the diff', 10), item('b-own', 'b-q', 'question', 'Which port?', 11));
    const side = await findRail();
    fireEvent.click(within(side).getByRole('link', { name: /Which port\?/ }));

    fireEvent.click(await within(side).findByRole('radio', { name: '8080' }));
    expect(within(side).queryByRole('textbox', { name: 'Message' })).toBeNull();
    expect(within(side).queryByRole('link', { name: 'Open bridge' })).toBeNull();
    // A shown ship turn would have asked for the conversation by now.
    expect(socket.sent.filter((m) => m.type === 'conversation_open')).toEqual([]);
  } finally {
    socket.stop();
  }
  fireEvent.click(within(rail()!).getByRole('button', { name: 'Send answers' }));

  const route = itemApi({ session: 'b-own' }, 'b-q', '/answer');
  await waitFor(() => expect(vi.mocked(api.call).mock.calls.filter(([method, path]) => method === 'POST' && path === route)).toHaveLength(1));
  await waitFor(() => expect(within(rail()!).getByRole('status').textContent).not.toBe(''));
  expect(waitingRow()).toBeNull();

  vi.useFakeTimers();
  const stop = watchAttention({ document: { title: '', querySelector: () => null }, navigator: {} });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(HOLD_MS + 1000);
  });
  stop();
  expect(rail()).toBeNull();
  expect(waitingRow()).not.toBeNull();
});

test('a ship with no Inbox items has no rail until it asks a question', async () => {
  board(shipOf('c-none', 'Quiet Seal'));
  expect(rail()).toBeNull();
  inboxItems.value = [item('c-none', 'c-none-q', 'question', 'Go on?', 10)];
  expect(await findRail()).toBeTruthy();
});

test('a review alone mounts no rail, and a question beside it does', async () => {
  const review = item('c-rev', 'c-rev-r', 'review', 'Review the diff', 10);
  board(shipOf('c-rev', 'Keen Tern'), review);
  expect(rail()).toBeNull();
  expect(waitingRow()).not.toBeNull();
  inboxItems.value = [review, item('c-rev', 'c-rev-q', 'question', 'Go on?', 11)];
  expect(await findRail()).toBeTruthy();
});

test('on a stacked layout a ship with an open question has no rail and says it waits on the Inbox', async () => {
  board(shipOf('c-narrow', 'Slim Gull'), item('c-narrow', 'c-narrow-q', 'question', 'Go on?', 10));
  await findRail();
  act(() => {
    media.stacked = true;
    media.listeners.forEach((fn) => fn());
  });
  await waitFor(() => expect(rail()).toBeNull());
  expect(waitingRow()).not.toBeNull();
});
