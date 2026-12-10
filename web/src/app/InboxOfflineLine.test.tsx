// A station's offline line reads from its facts in the viewer's zone, and one tap clears it.
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { clockTime } from './chat';
import type { Entry, InboxItem } from './inbox';
import { InboxPanel, Row } from './InboxPanel';
import { sharedInboxQueue } from './inbox';
import { go } from './router';
import { loadStation, thisStation } from './shipAddress';
import { inboxItems, inboxLoaded, offline, ships, shipsLoaded } from './shipsLink';
import { loadStations } from './stations';
import { surfaceById } from './surfaces';
import { STUDIO, stubStations, UNKNOWN } from './testStations';

// Local-zone times, so the clock the page shows is whatever zone the test runs in.
const NOW = new Date(2026, 11, 9, 15, 0);
const at = (d: number, h: number, m: number) => new Date(2026, 11, d, h, m);
const SINCE = at(9, 12, 2);
const BACK = at(9, 13, 10);
const EARLIER = at(5, 12, 2);
const remove = (id: string) => `/api/v1/inbox/_admiral/${id}/remove`;

type Facts = { since: Date; drops?: number; back?: Date };
const line = (id: string, f: Facts): InboxItem =>
  ({
    version: 1,
    id,
    session: '_admiral',
    kind: 'notice',
    created: f.since.toISOString(),
    title: 'SERVER TITLE',
    notice: { body: 'Went offline at 12:02 UTC', offline: { station: STUDIO, since: f.since.toISOString(), drops: f.drops ?? 1, ...(f.back ? { back: f.back.toISOString() } : {}) } },
  }) as unknown as InboxItem;

const entry = (id: string, f: Facts, over: Partial<Entry> = {}) =>
  ({ key: `item:_admiral/${id}`, type: 'item', session: '_admiral', id, folded: null, since: f.since.getTime(), item: line(id, f), ...over }) as unknown as Entry;

const row = (e: Entry, fold = vi.fn()) => render(<ul><Row e={e} now={NOW.getTime()} phone={false} selected={false} fold={fold} /></ul>);

beforeEach(async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(NOW);
  stubStations();
  await loadStation();
  await loadStations();
});
afterEach(() => {
  cleanup();
  // A folded row is held by the shared queue until its hold runs out, and the pinned clock never runs it out.
  sharedInboxQueue().tick(Infinity);
  go('/app/inbox', '');
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  inboxItems.value = [];
  inboxLoaded.value = false;
  offline.value = {};
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const text = () => screen.getByRole('listitem').textContent ?? '';
const stubRemove = (id: string, status = 200, body: unknown = {}) => {
  const sent: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (path: string, init: RequestInit = {}) => (sent.push(`${init.method ?? 'GET'} ${path}`), new Response(JSON.stringify(body), { status }))));
  return { sent, path: `POST ${remove(id)}` };
};

test('a station that dropped once reads "<name> went offline" from its facts, not the server title', () => {
  row(entry('offline-s-1', { since: SINCE }));
  expect(text()).toContain('Studio went offline');
  expect(text()).not.toContain('SERVER TITLE');
  expect(text()).not.toContain('times since');
});

test('a station that dropped again reads how many times since when it first went', () => {
  row(entry('offline-s-2', { since: SINCE, drops: 5 }));
  expect(text()).toContain(`Studio went offline · 5 times since ${clockTime(SINCE.toISOString())}`);
});

test('a station that came back reads the range it was away, with an en dash', () => {
  row(entry('offline-s-3', { since: SINCE, drops: 2, back: BACK }));
  expect(text()).toContain(`Studio was offline ${clockTime(SINCE.toISOString())}–${clockTime(BACK.toISOString())}`);
  expect(text()).not.toContain('went offline');
});

test('a drop on an earlier day names that day before the clock, in both the counted and the range forms', () => {
  const day = EARLIER.toLocaleDateString([], { month: 'short', day: 'numeric' });
  const clock = clockTime(EARLIER.toISOString());
  const { unmount } = row(entry('offline-s-4', { since: EARLIER, drops: 3 }));
  expect(text()).toMatch(new RegExp(`times since ${day}.*${clock}`));
  unmount();
  row(entry('offline-s-5', { since: EARLIER, back: BACK }));
  const backDay = BACK.toLocaleDateString([], { month: 'short', day: 'numeric' });
  expect(text()).toMatch(new RegExp(`was offline ${day}.*${clock}–${backDay}.*${clockTime(BACK.toISOString())}`));
});

test('a drop today carries no date', () => {
  row(entry('offline-s-6', { since: SINCE, drops: 2 }));
  expect(text()).toBe(`Studio went offline · 2 times since ${clockTime(SINCE.toISOString())}`);
});

test('the line is one button named for what a tap does, with nothing to expand', () => {
  row(entry('offline-s-7', { since: SINCE }));
  const b = screen.getByRole('button', { name: 'Clear: Studio went offline' });
  expect(b.hasAttribute('aria-expanded')).toBe(false);
  expect(screen.queryByRole('button', { name: 'Dismiss' })).toBeNull();
});

test('one tap sends one remove and folds the row, with no body to open first', async () => {
  const { sent, path } = stubRemove('offline-s-8');
  const fold = vi.fn();
  row(entry('offline-s-8', { since: SINCE }), fold);
  fireEvent.click(screen.getByRole('button', { name: /^Clear:/ }));
  await waitFor(() => expect(fold).toHaveBeenCalledWith('Removed from the inbox'));
  expect(sent).toEqual([path]);
  expect(screen.queryByText('Went offline at 12:02 UTC')).toBeNull();
});

test('a line the server will not remove shows why and stays', async () => {
  stubRemove('offline-s-9', 500, { error: 'disk is full' });
  const fold = vi.fn();
  row(entry('offline-s-9', { since: SINCE }), fold);
  fireEvent.click(screen.getByRole('button', { name: /^Clear:/ }));
  expect((await screen.findByRole('alert')).textContent).toBe('disk is full');
  expect(fold).not.toHaveBeenCalled();
});

const panel = async (items: InboxItem[], routes: Record<string, unknown> = {}) => {
  const server = stubStations(undefined, routes);
  vi.stubGlobal('WebSocket', class { readyState = 1; send() {} close() {} });
  await loadStations();
  inboxItems.value = items;
  inboxLoaded.value = true;
  shipsLoaded.value = true;
  go('/app/inbox', '');
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
  return server;
};

test('another drop updates the one row in place', async () => {
  await panel([line('offline-s-10', { since: SINCE })]);
  expect(screen.getAllByRole('button', { name: /^Clear:/ })).toHaveLength(1);
  await act(async () => {
    inboxItems.value = [line('offline-s-10', { since: SINCE, drops: 2 })];
  });
  const rows = screen.getAllByRole('button', { name: /^Clear:/ });
  expect(rows).toHaveLength(1);
  expect(rows[0].textContent).toContain(`2 times since ${clockTime(SINCE.toISOString())}`);
});

test('after a tap clears the line, the next drop shows as a new line at once', async () => {
  const server = await panel([line('offline-s-11', { since: SINCE })], { [remove('offline-s-11')]: {} });
  fireEvent.click(screen.getByRole('button', { name: /^Clear:/ }));
  await waitFor(() => expect(screen.getByRole('status').textContent).toBe('Removed from the inbox'));
  expect(server.sent).toContain(`POST ${remove('offline-s-11')}`);
  const again = at(9, 14, 30);
  await act(async () => {
    inboxItems.value = [line('offline-s-12', { since: again })];
  });
  expect(screen.getByRole('button', { name: 'Clear: Studio went offline' }).textContent).toContain('Studio went offline');
});

test('while its station is offline the line is live, not dimmed, and a tap still clears it', async () => {
  offline.value = { [STUDIO]: { seen: SINCE.toISOString() } };
  const server = await panel([line('offline-s-13', { since: SINCE })], { [remove('offline-s-13')]: {} });
  const b = screen.getByRole('button', { name: 'Clear: Studio went offline' });
  expect(b.getAttribute('aria-disabled')).toBeNull();
  expect(screen.getByRole('listitem').className).not.toMatch(/offline|dim|stale/);
  fireEvent.click(b);
  await waitFor(() => expect(screen.getByRole('status').textContent).toBe('Removed from the inbox'));
  expect(server.sent).toContain(`POST ${remove('offline-s-13')}`);
  expect(screen.getByRole('listitem').className).not.toMatch(/offline|dim|stale/);
});

test('a range that comes back on a later day names that day too', () => {
  const back = at(10, 9, 5);
  const now = at(10, 15, 0).getTime();
  const e = entry('offline-s-14', { since: at(9, 18, 0), back });
  render(<ul><Row e={e} now={now} phone={false} selected={false} fold={vi.fn()} /></ul>);
  const day = (d: Date) => d.toLocaleDateString([], { month: 'short', day: 'numeric' });
  expect(text()).toBe(`Studio was offline ${day(at(9, 18, 0))} ${clockTime(at(9, 18, 0).toISOString())}–${day(back)} ${clockTime(back.toISOString())}`);
});

test('an offline-shaped notice relayed from another station stays a plain notice', () => {
  row(entry('offline-s-15', { since: SINCE }, { station: STUDIO }));
  expect(screen.queryByRole('button', { name: /^Clear:/ })).toBeNull();
  expect(screen.getByRole('button').getAttribute('aria-expanded')).toBe('false');
});

test('a local notice with malformed offline facts stays a plain notice and does not throw', () => {
  for (const bad of [{ station: 1 }, 'x', true, { station: STUDIO, since: 5, drops: 1 }, { station: STUDIO, since: SINCE.toISOString(), drops: 'many' }, { station: STUDIO, since: SINCE.toISOString(), drops: 1, back: 7 }]) {
    const e = entry('offline-s-16', { since: SINCE });
    (e.item!.notice as { offline?: unknown }).offline = bad;
    const { unmount } = row(e);
    expect(screen.queryByRole('button', { name: /^Clear:/ })).toBeNull();
    unmount();
  }
});

test('while the remove is in flight the row shows it is busy, and a second tap sends nothing more', async () => {
  const sent: string[] = [];
  let release: (r: Response) => void = () => {};
  vi.stubGlobal('fetch', vi.fn((path: string, init: RequestInit = {}) => (sent.push(`${init.method ?? 'GET'} ${path}`), new Promise<Response>((r) => (release = r)))));
  row(entry('offline-s-17', { since: SINCE }));
  const b = screen.getByRole('button', { name: 'Clear: Studio went offline' });
  fireEvent.click(b);
  await waitFor(() => expect(b.getAttribute('aria-busy')).toBe('true'));
  expect(b.querySelector('.spinner')).not.toBeNull();
  fireEvent.click(b);
  expect(sent).toEqual([`POST ${remove('offline-s-17')}`]);
  await act(async () => release(new Response('{}', { status: 200 })));
});

test('an unpaired station reads by the name its facts carry, and with no name by its ID prefix', () => {
  const named = entry('offline-s-18', { since: SINCE });
  (named.item!.notice!.offline as { station: string; name?: string }).station = UNKNOWN;
  (named.item!.notice!.offline as { name?: string }).name = 'Old Laptop';
  const { unmount } = row(named);
  expect(text()).toBe('Old Laptop went offline');
  unmount();
  const bare = entry('offline-s-19', { since: SINCE });
  (bare.item!.notice!.offline as { station: string }).station = UNKNOWN;
  row(bare);
  expect(text()).toBe(`${UNKNOWN.slice(0, 6)} went offline`);
});

test('a paired station reads by its listed name, not the name in its facts', () => {
  const e = entry('offline-s-20', { since: SINCE });
  (e.item!.notice!.offline as { name?: string }).name = 'Stale Name';
  row(e);
  expect(text()).toBe('Studio went offline');
});

test('a facts name that is not a string makes the line plain', () => {
  const e = entry('offline-s-21', { since: SINCE });
  (e.item!.notice!.offline as { name?: unknown }).name = 7;
  row(e);
  expect(screen.queryByRole('button', { name: /^Clear:/ })).toBeNull();
});

// The server's push can take the item away before the remove's own response comes back.
const clearWithPushFirst = async (item: InboxItem, label: RegExp) => {
  await panel([item]);
  let release: (r: Response) => void = () => {};
  const real = globalThis.fetch;
  vi.stubGlobal('fetch', vi.fn((path: string, init?: RequestInit) => (String(path).endsWith('/remove') ? new Promise<Response>((r) => (release = r)) : real(path, init))));
  fireEvent.click(screen.getByRole('button', { name: label }));
  await act(async () => {
    inboxItems.value = [];
  });
  await act(async () => release(new Response('{}', { status: 200 })));
  await waitFor(() => expect(screen.getByRole('status').textContent).toBe('Removed from the inbox'));
};

test('a cleared line still shows the fold when the push that removes it lands before the response', async () => {
  await clearWithPushFirst(line('offline-s-22', { since: SINCE }), /^Clear:/);
});

test('a dismissed plain notice shows the fold when the push that removes it lands before the response', async () => {
  const plain = { ...line('plain-1', { since: SINCE }), notice: { body: 'Hello' }, title: 'Heads up' } as InboxItem;
  await panel([plain]);
  fireEvent.click(screen.getByRole('button', { name: /Heads up/ }));
  let release: (r: Response) => void = () => {};
  const real = globalThis.fetch;
  vi.stubGlobal('fetch', vi.fn((path: string, init?: RequestInit) => (String(path).endsWith('/remove') ? new Promise<Response>((r) => (release = r)) : real(path, init))));
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  await act(async () => {
    inboxItems.value = [];
  });
  await act(async () => release(new Response('{}', { status: 200 })));
  await waitFor(() => expect(screen.getByRole('status').textContent).toBe('Removed from the inbox'));
});
