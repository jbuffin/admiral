// An offline station's Inbox entries show dimmed, with answer and approve off and the reason shown.
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { HOLD_MS, sharedInboxQueue, type InboxItem } from './inbox';
import { InboxPanel } from './InboxPanel';
import { go, loc } from './router';
import { loadStation, thisStation } from './shipAddress';
import { chats, inboxItems, inboxLoaded, offline, ships, shipsLoaded, watchShips } from './shipsLink';
import { loadStations } from './stations';
import { surfaceById } from './surfaces';
import { SELF, ship, STUDIO, stubStations } from './testStations';

// Answers a conversation_open as the server does, so a Peek reads the page and a message box can appear.
class Socket {
  readyState = 1;
  onmessage?: (e: { data: string }) => void;
  send(data: string) {
    const { type, ship, station } = JSON.parse(data);
    if (type === 'conversation_open') queueMicrotask(() => this.onmessage?.({ data: JSON.stringify({ type: 'conversation_opened', ship, station }) }));
  }
  close() {}
}
let unwatch = () => {};

beforeEach(() => {
  offline.value = {};
});
afterEach(() => {
  cleanup();
  unwatch();
  // A folded row is held in the shared queue; let it expire so it doesn't count in the next test.
  sharedInboxQueue().tick(Date.now() + HOLD_MS + 1);
  go('/app/inbox', '');
  loc.value = { path: '/app/inbox', search: '' };
  offline.value = {};
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  inboxItems.value = [];
  inboxLoaded.value = false;
  chats.value = {};
  vi.unstubAllGlobals();
});

const REASON = 'Studio is offline';
const gone = { [STUDIO]: {} };
const relayed = `/api/v1/stations/${STUDIO}`;
const stale = { [STUDIO]: { name: 'Studio', missing: ['fleet-relay'] } };

async function open(path: string, list: Ship[], items: InboxItem[] = [], { phone = false, paired }: { phone?: boolean; paired?: Parameters<typeof stubStations>[0] } = {}) {
  const server = stubStations(paired);
  vi.stubGlobal('WebSocket', Socket);
  unwatch = watchShips();
  await loadStation();
  await loadStations();
  ships.value = list;
  shipsLoaded.value = true;
  inboxItems.value = items;
  inboxLoaded.value = true;
  go(path, '');
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={phone} />);
  return server;
}

const question = (session: string, id: string, name: string): InboxItem => ({
  version: 1,
  station: STUDIO,
  session,
  id,
  kind: 'question',
  created: '2026-11-01T10:00:00Z',
  title: 'Which port?',
  name,
  question: { questions: [{ id: 'p', text: 'Which port?', options: [{ label: '80' }, { label: '8080' }] }] },
});
const stop = (session: string, name: string, station = STUDIO) => ship(station, session, name, { status: 'needs_you', reason: 'stop', stop_since: '2026-11-01T10:00:00Z' });
const pr = { url: 'https://github.com/acme/api/pull/7', state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false, ready: true };
const mergeable = (session: string, name: string) => ship(STUDIO, session, name, { status: 'moored', stack_ready: true, merge_method: 'squash', prs: [pr] } as Partial<Ship>);

const rowOf = (name: RegExp) => screen.getByRole('link', { name }).closest('li')!;
const posts = (server: { sent: string[] }) => server.sent.filter((s) => s.startsWith('POST'));

test('an item row of an offline station is dimmed, and not once the station is online', async () => {
  offline.value = gone;
  await open('/app/inbox', [], [question('s-dim', 'q-dim', 'Gull')]);
  expect(rowOf(/Which port/).classList.contains('offline')).toBe(true);
  // The row stays listed and counted.
  expect(screen.getByRole('heading', { name: /Needs an answer/ }).textContent).toContain('1');
  act(() => {
    offline.value = {};
  });
  expect(rowOf(/Which port/).classList.contains('offline')).toBe(false);
});

test('a stop row of an offline station is dimmed, and its row still lists', async () => {
  offline.value = gone;
  await open('/app/inbox', [stop('s-dim-stop', 'Faraway')]);
  expect(rowOf(/Faraway/).classList.contains('offline')).toBe(true);
});

test('an online station’s rows are not dimmed beside an offline one’s', async () => {
  offline.value = gone;
  await open('/app/inbox', [stop('s-near', 'Nearby', SELF), stop('s-far', 'Faraway')]);
  expect(rowOf(/Nearby/).classList.contains('offline')).toBe(false);
  expect(rowOf(/Faraway/).classList.contains('offline')).toBe(true);
});

test('a merge row of an offline station is dimmed', async () => {
  offline.value = gone;
  await open('/app/inbox', [mergeable('s-merge-dim', 'Anchorage')]);
  expect(rowOf(/Anchorage/).classList.contains('offline')).toBe(true);
});

test('an offline station’s folded row is dimmed too', async () => {
  const path = `${relayed}/inbox/s-fold/q-fold/remove`;
  const server = stubStations(undefined, { [path]: {} });
  vi.stubGlobal('WebSocket', Socket);
  unwatch = watchShips();
  await loadStation();
  await loadStations();
  inboxItems.value = [question('s-fold', 'q-fold', 'Pelican')];
  inboxLoaded.value = true;
  shipsLoaded.value = true;
  go(`/app/stations/${STUDIO}/inbox/s-fold/item/q-fold`, '');
  render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Remove from inbox' }));
  fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
  await waitFor(() => expect(server.sent).toContain(`POST ${path}`));
  const folded = () => screen.queryAllByRole('status').map((s) => s.closest('li')!).find((li) => li.textContent?.includes('Pelican'));
  await waitFor(() => expect(folded()).toBeTruthy());
  expect(folded()!.classList.contains('offline')).toBe(false);
  act(() => {
    offline.value = gone;
  });
  expect(folded()!.classList.contains('offline')).toBe(true);
});

test('the phone list dims an offline station’s row', async () => {
  offline.value = gone;
  await open('/app/inbox', [], [question('s-phone', 'q-phone', 'Heron')], { phone: true });
  expect(rowOf(/Which port/).classList.contains('offline')).toBe(true);
});

test('an offline station’s question keeps Send answers and Remove from inbox off, and a tap says why', async () => {
  offline.value = gone;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-off/item/q-off`, [], [question('s-off', 'q-off', 'Gull')]);
  fireEvent.click(await screen.findByRole('radio', { name: '8080' }));
  const sendAnswers = screen.getByRole('button', { name: 'Send answers' });
  expect(sendAnswers.getAttribute('aria-disabled')).toBe('true');
  expect(screen.getByRole('button', { name: 'Remove from inbox' }).getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(sendAnswers);
  expect(screen.getByRole('tooltip').textContent).toBe(REASON);
  expect(posts(server)).toEqual([]);
});

test('a tap on Remove from inbox of an offline station says why and posts nothing', async () => {
  offline.value = gone;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-rm/item/q-rm`, [], [question('s-rm', 'q-rm', 'Gull')]);
  fireEvent.click(await screen.findByRole('button', { name: 'Remove from inbox' }));
  expect(screen.getByRole('tooltip').textContent).toBe(REASON);
  expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull();
  expect(posts(server)).toEqual([]);
});

test('offline outranks needs-an-update as the reason', async () => {
  offline.value = gone;
  await open(`/app/stations/${STUDIO}/inbox/s-both/item/q-both`, [], [question('s-both', 'q-both', 'Gull')], { paired: stale });
  fireEvent.click(await screen.findByRole('radio', { name: '8080' }));
  fireEvent.click(screen.getByRole('button', { name: 'Send answers' }));
  expect(screen.getByRole('tooltip').textContent).toBe(REASON);
});

test('an offline station’s Merge is off with the reason', async () => {
  offline.value = gone;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-merge/merge`, [mergeable('s-merge', 'Anchorage')]);
  const merge = await screen.findByRole('button', { name: 'Merge' });
  expect(merge.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(merge);
  expect(screen.getByRole('tooltip').textContent).toBe(REASON);
  expect(posts(server)).toEqual([]);
});

test('an offline station’s stop Peek says it is offline instead of opening the conversation', async () => {
  offline.value = gone;
  await open('/app/inbox', [stop('s-conv', 'Faraway')]);
  fireEvent.click(screen.getByRole('link', { name: /Faraway/ }));
  const peek = await screen.findByRole('region', { name: 'Peek' });
  expect(peek.textContent).toContain(REASON);
  expect(screen.queryByRole('textbox', { name: 'Message' })).toBeNull();
});

test('leaving an offline station’s stop sends no seen mark', async () => {
  offline.value = gone;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-quiet`, [stop('s-quiet', 'Faraway')]);
  await screen.findByRole('region', { name: 'Peek' });
  go('/app/inbox', '');
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Peek' })).toBeNull());
  expect(server.sent.filter((s) => s.endsWith('/seen'))).toEqual([]);
});

test('a question’s Peek re-enables its buttons when the station returns', async () => {
  offline.value = gone;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-back/item/q-back`, [], [question('s-back', 'q-back', 'Gull')]);
  fireEvent.click(await screen.findByRole('radio', { name: '8080' }));
  const peek = screen.getByRole('region', { name: 'Peek' });
  expect(screen.getByRole('button', { name: 'Send answers' }).getAttribute('aria-disabled')).toBe('true');
  act(() => {
    offline.value = {};
  });
  // The same Peek stays mounted: a return re-enables with no reload.
  expect(screen.getByRole('region', { name: 'Peek' })).toBe(peek);
  expect(screen.getByRole('button', { name: 'Send answers' }).getAttribute('aria-disabled')).not.toBe('true');
  expect(screen.getByRole('button', { name: 'Remove from inbox' }).getAttribute('aria-disabled')).not.toBe('true');
  expect(posts(server)).toEqual([]);
});

test('a stop Peek whose station returns shows the message box again', async () => {
  offline.value = gone;
  await open('/app/inbox', [stop('s-return', 'Faraway')]);
  fireEvent.click(screen.getByRole('link', { name: /Faraway/ }));
  await screen.findByRole('region', { name: 'Peek' });
  expect(screen.queryByRole('textbox', { name: 'Message' })).toBeNull();
  act(() => {
    offline.value = {};
  });
  expect(await screen.findByRole('textbox', { name: 'Message' })).toBeTruthy();
});

test('an offline question whose ship is still listed keeps its form, off with the reason, and opens no conversation', async () => {
  offline.value = gone;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-kept/item/q-kept`, [ship(STUDIO, 's-kept', 'Gull')], [question('s-kept', 'q-kept', 'Gull')]);
  fireEvent.click(await screen.findByRole('radio', { name: '8080' }));
  expect(screen.getByRole('region', { name: 'Peek' }).textContent).toContain(REASON);
  expect(screen.getByRole('button', { name: 'Send answers' }).getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(screen.getByRole('button', { name: 'Remove from inbox' }));
  expect(screen.getByRole('tooltip').textContent).toBe(REASON);
  expect(screen.queryByRole('textbox', { name: 'Message' })).toBeNull();
  go('/app/inbox', '');
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Peek' })).toBeNull());
  expect(posts(server)).toEqual([]);
});

test('the E key does not open the remove confirm of an offline station’s item', async () => {
  offline.value = gone;
  await open(`/app/stations/${STUDIO}/inbox/s-key/item/q-key`, [], [question('s-key', 'q-key', 'Gull')]);
  await screen.findByRole('button', { name: 'Remove from inbox' });
  fireEvent.keyDown(document.body, { key: 'e' });
  expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull();
});

test('leaving an offline station’s Ready to merge Peek sends no ready-seen mark', async () => {
  offline.value = gone;
  const server = await open(`/app/stations/${STUDIO}/inbox/s-rdy/merge`, [{ ...mergeable('s-rdy', 'Anchorage'), moored_at: '2026-11-01T10:00:00Z' } as Ship]);
  await screen.findByRole('button', { name: 'Merge' });
  go('/app/inbox', '');
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Peek' })).toBeNull());
  expect(server.sent.filter((s) => s.endsWith('/ready-seen'))).toEqual([]);
});

const notice = (session: string, id: string, station = STUDIO): InboxItem => ({ version: 1, station, session, id, kind: 'notice', created: '2026-11-01T10:00:00Z', title: 'Report saved', notice: { body: 'The report is in the repo.' } });
const openNotice = async () => {
  fireEvent.click(await screen.findByRole('button', { name: /Report saved/ }));
  return screen.getByRole('button', { name: 'Dismiss' });
};

test.each([
  ['is offline', REASON],
  ['needs an update', 'Studio needs an update for this'],
] as const)('the notice of a station that %s keeps Dismiss off, and a tap says why', async (state, said) => {
  if (state === 'is offline') offline.value = gone;
  const server = await open('/app/inbox', [], [notice('s-note', 'n-off')], { paired: state === 'is offline' ? undefined : stale });
  const dismiss = await openNotice();

  expect(dismiss.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(dismiss);
  expect(screen.getByRole('tooltip').textContent).toBe(said);
  expect(posts(server)).toEqual([]);
});

test.each([
  ['this station', SELF],
  ['a reachable, current station', STUDIO],
] as const)('the notice of %s keeps Dismiss on', async (state, station) => {
  if (state === 'this station') offline.value = gone;
  await open('/app/inbox', [], [notice('s-note', 'n-on', station)]);
  expect((await openNotice()).getAttribute('aria-disabled')).not.toBe('true');
});

test('the offline line about a station stays clearable while that station is offline', async () => {
  offline.value = gone;
  const line: InboxItem = { version: 1, station: SELF, session: '_admiral', id: 'offline-s-9', kind: 'notice', created: '2026-11-01T10:00:00Z', title: 'Studio went offline', notice: { body: 'Went offline at 10:00 UTC', offline: { station: STUDIO, since: '2026-11-01T10:00:00Z', drops: 1 } } };
  await open('/app/inbox', [], [line]);
  expect((await screen.findByRole('button', { name: /^Clear:/ })).getAttribute('aria-disabled')).not.toBe('true');
});
