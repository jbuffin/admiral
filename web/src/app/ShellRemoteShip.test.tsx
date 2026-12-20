// Boarding another station's ship: what the message box and the terminal send goes to that station.
import { act, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { InboxItem } from './inbox';
import type { MooredPR, PRDetail, Ship } from './api';
import { fleets, loaded } from './fleets';
import { go, loc } from './router';
import { Shell } from './Shell';
import { loadStation, thisStation } from './shipAddress';
import { inboxItems, inboxLoaded, ships, shipsFresh, shipsLoaded, watchShips } from './shipsLink';
import { loadStations } from './stations';
import { FakeSocket, SELF, ship, STUDIO, stubStations } from './testStations';

// xterm needs a real canvas; the sockets are what these tests look at.
vi.mock('../terminal', () => ({
  createTerminal: async () => ({ setStdin() {}, fit: () => undefined, dispose() {}, text: () => '', onData() {}, size: () => ({ cols: 80, rows: 24 }), join() {}, follow() {}, write() {}, focus() {} }),
}));

let stopShips: (() => void) | undefined;

beforeEach(() => {
  FakeSocket.all = [];
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [], limits: {}, sentences: [] } as never];
  loaded.value = true;
  vi.stubGlobal('WebSocket', FakeSocket);
});
afterEach(() => {
  stopShips?.();
  stopShips = undefined;
  vi.useRealTimers();
  thisStation.value = '';
  ships.value = [];
  inboxItems.value = [];
  inboxLoaded.value = false;
  shipsLoaded.value = false;
  shipsFresh.value = false;
  fleets.value = [];
  loaded.value = false;
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

const boat = { name: 'scout', conversation: true, harness: 'claude', status: 'underway', exit_code: null, exit_signal: null, launched: '2026-11-01T10:00:00Z' };
const twins = (session: string, faraway: Partial<Ship> = {}): Ship[] => [
  ship(SELF, session, 'Nearby', { crew: [boat], crew_live: 1 }),
  ship(STUDIO, session, 'Faraway', { crew: [boat], crew_live: 1, ...faraway }),
];

// The station list is this test's own, so a session's skills are never answered from another test's cache.
async function board(session: string, crew?: string, search = '', { faraway = {} as Partial<Ship>, routes = {} as Record<string, unknown> } = {}) {
  const at = `/api/v1/stations/${STUDIO}/ships/${session}${crew ? `/crew/${crew}` : ''}`;
  const server = stubStations(undefined, {
    // A terminal's reconnect check asks the opened station, which must answer.
    '/api/v1/ships': { ships: [] },
    [`${at}/conversation`]: { state: 'ok', items: [], more: false },
    [`${at}/messages`]: {},
    [`${at}/interrupt`]: {},
    [`${at}/skills`]: { mark: '/', skills: [{ name: 'tdd', description: 'Test first' }] },
    [`${at}/stop`]: {},
    [`${at}/return`]: {},
    [`${at}/wake`]: {},
    ...routes,
  });
  await loadStation();
  await loadStations();
  stopShips = watchShips();
  const socket = FakeSocket.ships()[0];
  socket.onopen?.();
  ships.value = twins(session, faraway);
  shipsLoaded.value = true;
  shipsFresh.value = true;
  go(`/app/stations/${STUDIO}/ships/${session}`, `?fleet=zulu${search}`);
  render(<Shell />);
  await screen.findByRole('tablist', { name: 'Faraway views' });
  if (crew) fireEvent.click(within(screen.getByRole('radiogroup', { name: 'Flotilla' })).getByRole('radio', { name: new RegExp(crew) }));
  const named = crew ? { crew } : {};
  const acknowledge = async () => {
    await vi.waitFor(() => expect(socket.sent).toContainEqual({ type: 'conversation_open', ship: session, station: STUDIO, ...named }));
    act(() => socket.receive({ type: 'conversation_opened', ship: session, station: STUDIO, ...named }));
    await vi.waitFor(() => expect(server.sent).toContain(`GET ${at}/conversation`));
  };
  const type = (text: string) => fireEvent.input(screen.getByRole('textbox', { name: 'Message' }), { target: { value: text } });
  // The same-named ship here must get none of it.
  const local = () => server.sent.filter((r) => new RegExp(`/api(/v1)?/(ships|inbox)/${session}(/|$)`).test(r));
  return { server, socket, at, acknowledge, type, local };
}

test.each([
  ['ship', 'm-1', undefined],
  ['crew boat', 'm-2', 'scout'],
])('a message, an interrupt and the skill list for a remote %s go to its station', async (_, session, crew) => {
  const { server, at, acknowledge, type, local } = await board(session, crew);
  await acknowledge();

  type('/');
  await screen.findByRole('listbox', { name: 'Skills' });
  expect(server.sent).toContain(`GET ${at}/skills`);

  type('hold fast');
  fireEvent.click(screen.getByRole('button', { name: 'Send' }));
  await vi.waitFor(() => expect(server.sent).toContain(`POST ${at}/messages`));

  const interrupt = screen.getByRole('button', { name: 'Interrupt' }) as HTMLButtonElement;
  await vi.waitFor(() => expect(interrupt.disabled).toBe(false));
  fireEvent.click(interrupt);
  await vi.waitFor(() => expect(server.sent).toContain(`POST ${at}/interrupt`));
  expect(local()).toEqual([]);
});

test.each([
  ['a picked crew boat', 'p-1', 'scout', true],
  ['the ship itself', 'p-2', undefined, false],
])('whether %s has an access strip above its conversation', async (_, session, crew, shown) => {
  await board(session, crew);
  expect(screen.queryByText(/on Claude ·/) !== null).toBe(shown);
});

test('every request for a boarded remote ship goes under its station', async () => {
  const { server, acknowledge, local } = await board('m-3');
  await acknowledge();
  const under = `/api/v1/stations/${STUDIO}/ships/m-3`;
  await vi.waitFor(() => expect(server.sent).toContain(`GET ${under}/usage`));
  fireEvent.click(screen.getByRole('tab', { name: /^Agents/ }));
  await new Promise((r) => setTimeout(r));
  expect(server.sent.filter((r) => r.includes('/m-3') && !r.split(' ')[1].startsWith(`${under}/`))).toEqual([]);
  expect(local()).toEqual([]);
});

test.each([
  ['ship', 't-1', undefined, ''],
  ['crew boat', 't-2', 'scout', '/crew/scout'],
])('the terminal of a remote %s joins through the opened station and rejoins after a drop', async (_, session, crew, under) => {
  await board(session, crew, '&tab=terminal');
  if (crew) fireEvent.click(screen.getByRole('tab', { name: 'Terminal' }));
  const path = `/ws/v1/stations/${STUDIO}/bridge/${session}${under}`;
  const joined = () => FakeSocket.bridges().filter((s) => new URL(s.url).pathname === path);
  await vi.waitFor(() => expect(joined()).toHaveLength(1));
  vi.useFakeTimers();
  act(() => joined()[0].drop());
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1000);
  });
  expect(joined()).toHaveLength(2);
  expect(FakeSocket.bridges().filter((s) => new URL(s.url).pathname.startsWith('/ws/v1/bridge/'))).toEqual([]);
});

const button = (name: string) => screen.getByRole('button', { name });
const confirm = async (sheet: string, choice = sheet) => fireEvent.click(within(await screen.findByRole('dialog', { name: sheet })).getByRole('button', { name: choice }));
const under = (session: string) => `/api/v1/stations/${STUDIO}/ships/${session}`;

test("another station's ship offers Return to port, Hand to Commodore and Stop ship, and no Open in VS Code", async () => {
  await board('a-1', undefined, '', { faraway: { dir: '/Users/far/repo' } });
  for (const name of ['Return to port', 'Hand to Commodore', 'Stop ship']) expect(button(name)).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Open in VS Code' })).toBeNull();
});

test.each([
  ['Stop ship', 'a-2', 'stop'],
  ['Return to port', 'a-3', 'return'],
])("%s on another station's ship goes to its station once confirmed", async (name, session, action) => {
  const { server, local } = await board(session);
  fireEvent.click(button(name));
  await confirm(name);
  await vi.waitFor(() => expect(server.sent).toContain(`POST ${under(session)}/${action}`));
  expect(local()).toEqual([]);
});

test("another station's ship with open PRs is offered Moor from the stop sheet, at its station", async () => {
  const { server, local } = await board('a-4', undefined, '', { faraway: { open_prs: ['https://github.com/acme/api/pull/7'] } });
  fireEvent.click(button('Stop ship'));
  await confirm('Stop ship', 'Moor');
  await vi.waitFor(() => expect(server.sent).toContain(`POST ${under('a-4')}/stop`));
  expect(local()).toEqual([]);
});

test("another station's moored ship is woken at its station", async () => {
  const { server, local } = await board('a-5', undefined, '', { faraway: { status: 'moored' } });
  fireEvent.click(button('Wake'));
  await vi.waitFor(() => expect(server.sent).toContain(`POST ${under('a-5')}/wake`));
  expect(local()).toEqual([]);
});

test("a Stop the ship's station can't be reached for says so in the sheet and leaves the ship up", async () => {
  const offline = new Response(JSON.stringify({ error: 'Studio is offline' }), { status: 502 });
  await board('a-6', undefined, '', { routes: { [`${under('a-6')}/stop`]: offline } });
  fireEvent.click(button('Stop ship'));
  await confirm('Stop ship');
  const sheet = screen.getByRole('dialog', { name: 'Stop ship' });
  expect((await within(sheet).findByRole('alert')).textContent).toBe('Studio is offline');
  expect(loc.value.path).toBe(`/app/stations/${STUDIO}/ships/a-6`);
  expect(screen.getByRole('tablist', { name: 'Faraway views' })).toBeTruthy();
});

test("on the phone another station's ship has Stop ship in its More actions menu", async () => {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 640px)', addEventListener() {}, removeEventListener() {} }));
  const { server } = await board('a-7');
  fireEvent.click(button('More actions'));
  fireEvent.click(screen.getByRole('menuitem', { name: 'Stop ship' }));
  await confirm('Stop ship');
  await vi.waitFor(() => expect(server.sent).toContain(`POST ${under('a-7')}/stop`));
});

const PR_URL = 'https://github.com/acme/api/pull/7';
const readyPR: MooredPR = { url: PR_URL, state: 'OPEN', review: 'APPROVED', checks: 'SUCCESS', mergeable: 'MERGEABLE', conflicts: false, behind: false, ready: true, merge_reasons: [] } as MooredPR;
const prDetail = { number: 7, url: PR_URL, title: 'Add the far thing', body: '', state: 'OPEN', draft: false, head: 'thing', base: 'main', review: 'APPROVED', checks: 'SUCCESS', mergeable: 'MERGEABLE', merge_state: 'CLEAN', failing_checks: [], reviews: [], requested: [], threads: [], comments: [], stack: null } as unknown as PRDetail;

test("another station's ship with an open PR has the PR tab and a PR summary in its header, and the tab reads that station's PR", async () => {
  const { server, local } = await board('pr-1', undefined, '', { faraway: { prs: [readyPR] }, routes: { [`${under('pr-1')}/pr`]: prDetail } });
  expect(await screen.findByText(/Ready to merge/)).toBeTruthy();
  fireEvent.click(screen.getByRole('tab', { name: /^PR/ }));
  expect(await screen.findByText('Add the far thing')).toBeTruthy();
  expect(server.sent).toContain(`GET ${under('pr-1')}/pr`);
  expect(local()).toEqual([]);
});

const waiting = (session: string, kind: 'question' | 'review', title: string) =>
  ({
    id: `${session}-i`,
    station: STUDIO,
    session,
    name: 'Faraway',
    kind,
    title,
    version: 1,
    created: '2026-01-01T09:00:00Z',
    ...(kind === 'question' ? { question: { questions: [{ id: 'p', text: title, options: [{ label: 'Yes' }] }] } } : { review: { summary: title } }),
  }) as unknown as InboxItem;

test("another station's ship with an open Inbox item shows the cue above its message box", async () => {
  await board('ib-1');
  inboxItems.value = [waiting('ib-1', 'review', 'Look at the far diff')];
  inboxLoaded.value = true;
  expect(await screen.findByText('Waiting on the Inbox')).toBeTruthy();
  expect(screen.getByText(/Look at the far diff/)).toBeTruthy();
  const go = screen.getByRole('link', { name: 'Go to Inbox' });
  expect(go.getAttribute('href')).toMatch(new RegExp(`^/app/stations/${STUDIO}/inbox/ib-1/item/`));
});

test("another station's ship with an open question shows it in the ship's Inbox rail, and a same-session item of this station's is not there", async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  await board('ib-2');
  const here = { ...waiting('ib-2', 'question', 'A question for here'), station: SELF, id: 'ib-2-here' };
  inboxItems.value = [waiting('ib-2', 'question', 'A question out there'), here];
  inboxLoaded.value = true;
  const rail = (await screen.findByText(/^Inbox · Faraway/)).closest('aside') as HTMLElement;
  expect(within(rail).getByText(/A question out there/)).toBeTruthy();
  expect(within(rail).queryByText(/A question for here/)).toBeNull();
});
