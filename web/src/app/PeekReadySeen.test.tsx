// Leaving Peek on a "Ready to merge" entry tells the server it has been seen; leaving any other Peek does not.
import { cleanup, render, waitFor } from '@testing-library/preact';
import { render as renderUnflushed } from 'preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import type { Entry } from './inbox';
import { Peek } from './Peek';
import { loc } from './router';
import { ships } from './shipsLink';

const start = ships.value;
const startLoc = loc.value;
let posts: { path: string; body: unknown }[] = [];
beforeEach(() => {
  posts = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      if (init?.method === 'POST') posts.push({ path, body: init.body ? JSON.parse(init.body as string) : undefined });
      return new Response(JSON.stringify({ shape: 'single', prs: [] }));
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  ships.value = start;
  loc.value = startLoc;
});

const MOORED_AT = '2026-12-01T10:00:00Z';
const shipOf = (session: string, extra: Record<string, unknown> = {}) =>
  ({ session, name: session, status: 'moored', stack_ready: true, moored_at: MOORED_AT, merge_method: 'squash', crew: [], prs: [{ url: 'https://github.com/o/api/pull/7' }], ...extra }) as unknown as Ship;
const mergeEntry = (ship: Ship) => ({ key: `merge:${ship.session}`, type: 'merge', session: ship.session, ship, folded: null, since: 0 }) as unknown as Entry;

function open(entry: Entry) {
  return render(<Peek entry={entry} fold={vi.fn()} />);
}

// Outside act, so the leave lands before Preact has run any passive effect, as a quick tap on Back does.
function openAndLeaveAtOnce(entry: Entry) {
  const root = document.createElement('div');
  renderUnflushed(<Peek entry={entry} fold={vi.fn()} />, root);
  renderUnflushed(null, root);
}

const readySeen = () => posts.filter((p) => p.path.endsWith('/ready-seen'));

/** Leaves a Peek that must post, so a Peek left before it has had the same chance to. */
async function leaveAReadyEntry(session: string) {
  const ship = shipOf(session);
  ships.value = [...ships.value, ship];
  open(mergeEntry(ship)).unmount();
  await waitFor(() => expect(readySeen().map((p) => p.path)).toContain(`/api/v1/ships/${session}/ready-seen`));
}

test('leaving Peek on a ready entry posts ready-seen once with the mooring it showed', async () => {
  const ship = shipOf('calm-otter');
  ships.value = [ship];
  const peek = open(mergeEntry(ship));
  expect(readySeen()).toEqual([]);

  peek.unmount();
  await waitFor(() => expect(readySeen()).toEqual([{ path: '/api/v1/ships/calm-otter/ready-seen', body: { moored_at: MOORED_AT } }]));
});

test.each([
  ['stopped being ready', { stack_ready: false }],
  ['was already seen', { ready_seen: true }],
  ['moored again', { moored_at: '2026-12-01T11:00:00Z' }],
])('a ship that %s while Peek was open is not marked on leaving', async (_, change) => {
  const ship = shipOf('calm-otter');
  ships.value = [ship];
  const peek = open(mergeEntry(ship));
  ships.value = [shipOf('calm-otter', change)];
  peek.unmount();

  await leaveAReadyEntry('witness');
  expect(readySeen().filter((p) => p.path.includes('calm-otter'))).toEqual([]);
});

test('leaving Peek on a question of a ready ship does not mark its ready entry', async () => {
  ships.value = [shipOf('calm-otter')];
  const question = { key: 'item:calm-otter/q-1', type: 'item', session: 'calm-otter', id: 'q-1', folded: null, since: 0, item: { id: 'q-1', session: 'calm-otter', kind: 'question', name: 'calm-otter', title: 'Which port?', question: { questions: [] } } } as unknown as Entry;
  open(question).unmount();

  await leaveAReadyEntry('witness');
  expect(readySeen().filter((p) => p.path.includes('calm-otter'))).toEqual([]);
});

test('leaving Peek on a stop marks the stop seen and not any ready entry', async () => {
  const ship = shipOf('calm-otter', { status: 'needs_you', reason: 'question', stop_since: MOORED_AT, stack_ready: true });
  ships.value = [ship];
  open({ key: 'stop:calm-otter', type: 'stop', session: 'calm-otter', ship, folded: null, since: 0 } as unknown as Entry).unmount();
  await waitFor(() => expect(posts.map((p) => p.path)).toContain('/api/v1/ships/calm-otter/seen'));

  await leaveAReadyEntry('witness');
  expect(readySeen().filter((p) => p.path.includes('calm-otter'))).toEqual([]);
});

test('a Peek remounted while the path still names the entry marks nothing', async () => {
  const ship = shipOf('calm-otter');
  ships.value = [ship];
  loc.value = { path: '/app/inbox/calm-otter/merge', search: '' };
  open(mergeEntry(ship)).unmount();

  await leaveAReadyEntry('witness');
  expect(readySeen().filter((p) => p.path.includes('calm-otter'))).toEqual([]);
});

test.each([
  ['ready entry', 'ready-seen', {}, 'merge'],
  ['stop', 'seen', { status: 'needs_you', reason: 'question', stop_since: MOORED_AT }, 'stop'],
])('a %s left as soon as Peek opens is still marked', async (_, route, change, type) => {
  const ship = shipOf('calm-otter', change);
  ships.value = [ship];
  openAndLeaveAtOnce({ ...mergeEntry(ship), key: `${type}:calm-otter`, type } as Entry);

  await waitFor(() => expect(posts.map((p) => p.path)).toContain(`/api/v1/ships/calm-otter/${route}`));
});
