/** The Inbox entry for lost ships: its words, its list, each ship's action and Resume all. */
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { InboxPanel } from './InboxPanel';
import { go } from './router';
import { loadStation, thisStation } from './shipAddress';
import { inboxItems, inboxLoaded, offline, ships, shipsLoaded, watchShips } from './shipsLink';
import { loadStations } from './stations';
import { surfaceById } from './surfaces';
import { FakeSocket, SELF, ship, STUDIO } from './testStations';

let unwatch = () => {};

afterEach(() => {
  cleanup();
  unwatch();
  go('/app/inbox', '');
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  offline.value = {};
  inboxItems.value = [];
  inboxLoaded.value = false;
  vi.unstubAllGlobals();
});

const lost = (session: string, name: string, recover?: 'resume' | 'fresh', station = SELF) =>
  ship(station, session, name, { status: 'lost', lost_at: '2026-12-01T10:00:00Z', recover });

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
type Answer = (path: string) => Response | Promise<Response>;

const mount = () => render(<InboxPanel surface={surfaceById('inbox')} title={false} phone={false} />);

async function open(list: Ship[], answer: Answer = () => json({}, 201)) {
  const posts: string[] = [];
  const self = { id: SELF, name: 'MacBook Pro' };
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    const path = new URL(url, 'http://admiral.test').pathname;
    if (init.method === 'POST') {
      if (/\/(resume|relaunch|dismiss)$/.test(path)) posts.push(path);
      return answer(path);
    }
    if (path === '/api/v1/version') return json({ station: self });
    if (path === '/api/v1/stations') return json({ self, stations: [{ id: STUDIO, name: 'Studio' }] });
    return json({}, 404);
  });
  unwatch = watchShips();
  await loadStation();
  await loadStations();
  ships.value = list;
  shipsLoaded.value = true;
  inboxLoaded.value = true;
  go('/app/inbox', '');
  mount();
  return posts;
}

const openEntry = (name = /ships? (was|were) lost/) => {
  fireEvent.click(screen.getByRole('link', { name }));
  return screen.getByRole('region', { name: 'Peek' });
};
const rowOf = (peek: HTMLElement, name: string) => {
  const row = within(peek).getAllByRole('listitem').find((li) => li.textContent?.includes(name));
  expect(row, `the list has ${name}`).toBeTruthy();
  return within(row!);
};
const resumeAll = () => screen.queryByRole('button', { name: 'Resume all' });

test.each([
  ['one lost ship', [lost('s-a', 'Able', 'resume')], /1 ship was lost/],
  ['two lost ships', [lost('s-a', 'Able', 'resume'), lost('s-b', 'Baker', 'fresh')], /2 ships were lost/],
])('%s: one entry that needs an answer', async (_, list, words) => {
  await open(list);
  expect(screen.getByRole('link', { name: words })).toBeTruthy();
  const answer = screen.getByRole('region', { name: /Needs an answer/ });
  expect(within(answer).getAllByRole('link')).toHaveLength(1);
  expect(within(answer).getByRole('link', { name: words })).toBeTruthy();
});

test('the entry lists each lost ship with its own action and Dismiss', async () => {
  await open([lost('s-a', 'Able', 'resume'), lost('s-b', 'Baker', 'fresh'), lost('s-c', 'Cable')]);
  const peek = openEntry();
  const offered = (name: string) => ['Resume', 'Relaunch fresh', 'Dismiss'].filter((n) => rowOf(peek, name).queryByRole('button', { name: n }));
  expect(offered('Able')).toEqual(['Resume', 'Dismiss']);
  expect(offered('Baker')).toEqual(['Relaunch fresh', 'Dismiss']);
  expect(offered('Cable')).toEqual(['Dismiss']);
});

test('the list says on a ship’s own row that bringing it back failed', async () => {
  await open([lost('s-a', 'Able', 'resume'), { ...lost('s-b', 'Baker', 'fresh'), resume_failed: true, failed_exit: 3 }]);
  const peek = openEntry();
  const failed = /harness exited before the conversation started \(exit code 3\)/;
  expect(rowOf(peek, 'Baker').getByText(failed)).toBeTruthy();
  expect(rowOf(peek, 'Able').queryByText(failed)).toBeNull();
});

test('a ship resumed from the list posts for that ship only', async () => {
  const posts = await open([lost('s-a', 'Able', 'resume'), lost('s-b', 'Baker', 'resume')]);
  fireEvent.click(rowOf(openEntry(), 'Baker').getByRole('button', { name: 'Resume' }));
  await waitFor(() => expect(posts).toEqual(['/api/v1/ships/s-b/resume']));
});

test('Dismiss from the list asks first', async () => {
  const posts = await open([lost('s-a', 'Able')]);
  fireEvent.click(rowOf(openEntry(), 'Able').getByRole('button', { name: 'Dismiss' }));
  const sheet = await screen.findByRole('dialog');
  expect(sheet.textContent).toContain('Able');
  expect(posts).toEqual([]);
  fireEvent.click(within(sheet).getByRole('button', { name: 'Dismiss' }));
  await waitFor(() => expect(posts).toEqual(['/api/v1/ships/s-a/dismiss']));
});

test.each([
  ['some can resume', 'resume' as const, 'fresh' as const, true],
  ['all can only start fresh', 'fresh' as const, 'fresh' as const, false],
  ['none has an offer', undefined, undefined, false],
])('Resume all is offered only when %s', async (_, a, b, want) => {
  await open([lost('s-a', 'Able', a), lost('s-b', 'Baker', b)]);
  rowOf(openEntry(), 'Able');
  expect(resumeAll() !== null).toBe(want);
});

test('Resume all shows which ship did not come back and why, for as long as it is lost', async () => {
  const words = 'the folder of Baker is gone';
  const baker = lost('s-b', 'Baker', 'resume');
  const posts = await open([lost('s-a', 'Able', 'resume'), baker], () =>
    json({ ships: [{ session: 's-a', name: 'Able', ship: {} }, { session: 's-b', name: 'Baker', error: words }] }),
  );
  openEntry();
  fireEvent.click(screen.getByRole('button', { name: 'Resume all' }));
  await waitFor(() => expect(posts).toEqual(['/api/v1/lost/resume']));
  await waitFor(() => expect(screen.getByRole('region', { name: 'Peek' }).textContent).toContain(words));
  await act(async () => void (ships.value = [ship(SELF, 's-a', 'Able'), baker]));
  go('/app/inbox', '');
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Peek' })).toBeNull());
  expect(openEntry(/1 ship was lost/).textContent).toContain(words);
});

test('another station’s lost ships have an entry of their own that names it', async () => {
  await open([lost('s-a', 'Able', 'resume'), lost('s-f', 'Faraway', 'resume', STUDIO), lost('s-g', 'Gull', 'fresh', STUDIO)]);
  expect(screen.getByRole('link', { name: /1 ship was lost/ })).toBeTruthy();
  const away = screen.getByRole('link', { name: /2 ships were lost/ });
  expect(away.textContent).toContain('Studio');
  const href = away.getAttribute('href')!;
  cleanup();
  go(href, '');
  mount();
  const peek = screen.getByRole('region', { name: 'Peek' });
  rowOf(peek, 'Faraway');
  rowOf(peek, 'Gull');
  expect(peek.textContent).not.toContain('Able');
});

test('Resume all for another station resumes its ships one at a time and carries on past a failure', async () => {
  let release = (_: Response) => {};
  let calls = 0;
  const posts = await open(
    [lost('s-f', 'Faraway', 'resume', STUDIO), lost('s-g', 'Gull', 'fresh', STUDIO), lost('s-h', 'Heron', 'resume', STUDIO)],
    () => (++calls === 1 ? new Promise<Response>((r) => (release = r)) : json({}, 201)),
  );
  openEntry(/3 ships were lost/);
  fireEvent.click(screen.getByRole('button', { name: 'Resume all' }));
  await waitFor(() => expect(posts).toHaveLength(1));
  // Anything sent alongside the first would be out by now.
  await act(async () => {});
  expect(posts).toHaveLength(1);
  await act(async () => release(json({ error: 'that folder is gone' }, 409)));
  await waitFor(() => expect(posts).toHaveLength(2));
  expect([...posts].sort()).toEqual(['s-f', 's-h'].map((s) => `/api/v1/stations/${STUDIO}/ships/${s}/resume`));
  await waitFor(() => expect(screen.getByRole('region', { name: 'Peek' }).textContent).toContain('that folder is gone'));
});

test('an offline station has no lost entry', async () => {
  await open([lost('s-f', 'Faraway', 'resume', STUDIO)]);
  expect(screen.getByRole('link', { name: /1 ship was lost/ })).toBeTruthy();
  await act(async () => void (offline.value = { [STUDIO]: {} }));
  expect(screen.queryByRole('link', { name: /ships? (was|were) lost/ })).toBeNull();
});
