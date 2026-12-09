// The shell loads station names, and a ship's route shows its station and offers only what that station can do from here.
import { render, screen, within } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { fleets, loaded } from './fleets';
import { go, loc } from './router';
import { Shell } from './Shell';
import { loadStation, thisStation } from './shipAddress';
import { inboxItems, inboxLoaded, ships, shipsLoaded, watchShips } from './shipsLink';
import { loadStations } from './stations';
import { FakeSocket, SELF, ship, STUDIO, stubStations } from './testStations';

let stopShips: (() => void) | undefined;

beforeEach(() => {
  FakeSocket.all = [];
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [], limits: {}, sentences: [] } as never];
  loaded.value = true;
});
afterEach(() => {
  stopShips?.();
  stopShips = undefined;
  inboxItems.value = [];
  inboxLoaded.value = false;
  thisStation.value = '';
  ships.value = [];
  shipsLoaded.value = false;
  fleets.value = [];
  loaded.value = false;
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

const load = async () => {
  await loadStation();
  await loadStations();
};
const show = (path: string, list: Ship[]) => {
  ships.value = list;
  shipsLoaded.value = true;
  go(path, '?fleet=zulu');
  return render(<Shell />);
};
const header = (name: string) => screen.getByRole('heading', { name: new RegExp(`^${name}`) }).parentElement!;
const naming = (sent: string[], session: string) => sent.filter((r) => new RegExp(`/api(/v1)?(/stations/[0-9a-f]{32})?/ships/${session}(/|$)`).test(r));
const phone = () => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 640px)', addEventListener() {}, removeEventListener() {} }));
// Wide enough for the Inbox rail, which a stacked layout hides.
const wide = () => vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
const boarded = (name: string) => screen.findByRole('tablist', { name: `${name} views` });
const tabs = (list: HTMLElement) => within(list).getAllByRole('tab').map((t) => t.textContent);
const main = () => screen.getByRole('main');
const pr = { url: 'https://github.com/o/r/pull/7', state: 'OPEN', ready: true };
// Everything a live ship can offer, so a local one shows all of it and a remote one has something to hide.
const offering = { dir: '/Users/me/repo', prs: [pr], open_prs: [pr.url], hand_refusal: 'Finish the plan first.', hand_failed: 'the harness was busy' } as unknown as Partial<Ship>;
const editors = { '/api/v1/editors': { local: false, vscode: { installed: true } } };
const question = (station: string | undefined, session: string) =>
  ({ station, session, id: `q-${session}`, name: session, kind: 'question', title: 'Which port?', version: 1, created: '2026-11-01T10:00:00Z', question: { questions: [{ id: 'p', text: 'Which port?', options: [{ label: '80' }] }] } }) as never;
const HAND_NOTES = /Finish the plan first\.|Not handed to Commodore/;

test('the shell loads the station list when it starts, and again for a ship from a station not in it', async () => {
  const server = stubStations({});
  await loadStation();
  show('/app/ships', [ship(SELF, 's-1', 'Nearby')]);
  const loads = () => server.sent.filter((r) => r === 'GET /api/v1/stations').length;
  await vi.waitFor(() => expect(loads()).toBeGreaterThan(0));
  const first = loads();
  server.paired = { [STUDIO]: 'Studio' };
  // A ship on another station shows in this fleet's list when this fleet launched it there.
  ships.value = [ship(SELF, 's-1', 'Nearby'), ship(STUDIO, 's-2', 'Faraway', { fleet: 'far', launching_station: SELF, launching_fleet: 'zulu' })];
  await vi.waitFor(() => expect(loads()).toBeGreaterThan(first));
  await vi.waitFor(() => expect(screen.getByText('Studio')).toBeTruthy());
  expect(screen.getByText('MacBook Pro')).toBeTruthy();
});

test('a local route finds this station’s ship, not a remote one of the same session, and its flotilla names no station', async () => {
  stubStations();
  await load();
  const boat = { name: 'scout', conversation: true, harness: 'claude', status: 'underway', exit_code: null, exit_signal: null, launched: '2026-11-01T10:00:00Z' };
  show('/app/ships/s-1', [ship(STUDIO, 's-1', 'Faraway'), ship(SELF, 's-1', 'Nearby', { crew: [boat], crew_live: 1 })]);
  expect(within(header('Nearby')).getByText('MacBook Pro')).toBeTruthy();
  const flotilla = screen.getByRole('radiogroup', { name: 'Flotilla' });
  expect(flotilla.textContent).not.toContain('MacBook Pro');
  expect(screen.queryByRole('heading', { name: /Faraway/ })).toBeNull();
});

test('a ship with no station is this station’s', async () => {
  stubStations();
  await load();
  show('/app/ships/s-1', [ship(STUDIO, 's-1', 'Faraway'), ship(undefined, 's-1', 'Nearby')]);
  expect(screen.getByRole('heading', { name: /^Nearby/ })).toBeTruthy();
});

test('a local ship offers what the remote one below leaves out', async () => {
  wide();
  stubStations(undefined, editors);
  await load();
  inboxItems.value = [question(undefined, 'l-1')];
  inboxLoaded.value = true;
  show('/app/ships/l-1', [ship(SELF, 'l-1', 'Nearby', offering)]);
  expect(tabs(await boarded('Nearby'))).toEqual(['Conversation', 'Terminal', 'PR1', 'Agents']);
  for (const name of ['Return to port', 'Hand to Commodore', 'Open in VS Code', 'Stop ship']) expect(within(main()).getByRole('button', { name })).toBeTruthy();
  expect(within(main()).getByRole('button', { name: /View PRs/ })).toBeTruthy();
  expect(main().textContent).toMatch(HAND_NOTES);
  await vi.waitFor(() => expect(main().textContent).toContain('Not available for remote users yet.'));
  expect(await screen.findByRole('complementary', { name: 'Inbox' })).toBeTruthy();
});

test('on a phone a local ship’s head has the More actions menu', async () => {
  phone();
  stubStations();
  await load();
  show('/app/ships/l-2', [ship(SELF, 'l-2', 'Nearby', offering)]);
  await boarded('Nearby');
  expect(screen.getByRole('button', { name: 'More actions' })).toBeTruthy();
});

test('a remote ship’s route shows the ship view with its station, without the PR tab or what only its station can do', async () => {
  wide();
  const server = stubStations(undefined, editors);
  await load();
  // The inbox lists no remote items today; one here shows the rail and the cue are not rendered at all.
  inboxItems.value = [question(STUDIO, 'r-1')];
  inboxLoaded.value = true;
  show(`/app/stations/${STUDIO}/ships/r-1`, [ship(STUDIO, 'r-1', 'Faraway', offering)]);
  expect(tabs(await boarded('Faraway'))).toEqual(['Conversation', 'Terminal', 'Agents']);
  expect(within(main()).getByRole('textbox', { name: 'Message' })).toBeTruthy();
  expect(within(header('Faraway')).getByText('Studio')).toBeTruthy();
  await new Promise((r) => setTimeout(r));
  expect(within(main()).queryByRole('button', { name: /Wake|Return to port|Stop ship|Hand to Commodore|Open in VS Code|View PRs/ })).toBeNull();
  expect(within(main()).queryByRole('link', { name: /Open in VS Code|Go to Inbox/ })).toBeNull();
  expect(main().textContent).not.toMatch(HAND_NOTES);
  expect(main().textContent).not.toContain('Not available for remote users yet.');
  expect(screen.queryByRole('complementary', { name: 'Inbox' })).toBeNull();
  expect(server.sent).not.toContain('GET /api/v1/editors');
});

test('a remote ship’s route asked to open on PR opens on Conversation', async () => {
  stubStations();
  await load();
  ships.value = [ship(STUDIO, 'r-2', 'Faraway', offering)];
  shipsLoaded.value = true;
  go(`/app/stations/${STUDIO}/ships/r-2`, '?fleet=zulu&tab=pr');
  render(<Shell />);
  const list = await boarded('Faraway');
  expect(within(list).getByRole('tab', { selected: true }).textContent).toBe('Conversation');
});

test('on a phone a remote ship’s head has no More actions menu', async () => {
  phone();
  stubStations();
  await load();
  show(`/app/stations/${STUDIO}/ships/r-3`, [ship(STUDIO, 'r-3', 'Faraway', offering)]);
  await boarded('Faraway');
  expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
});

test.each([
  ['with nothing recorded', []],
  ['with a conversation to show', [{ id: 'a1', kind: 'assistant', text: 'Opened the PR.', at: '2026-11-01T10:00:00Z' }]],
])('a moored remote ship %s says to wake it on its station and has no message box', async (_, items) => {
  const page = { state: items.length ? 'ok' : 'none', items, more: false };
  stubStations(undefined, { [`/api/v1/stations/${STUDIO}/ships/r-4/conversation`]: page });
  await load();
  vi.stubGlobal('WebSocket', FakeSocket);
  stopShips = watchShips();
  FakeSocket.ships()[0].onopen?.();
  show(`/app/stations/${STUDIO}/ships/r-4`, [ship(STUDIO, 'r-4', 'Faraway', { status: 'moored', stack_ready: true })]);
  await boarded('Faraway');
  FakeSocket.ships()[0].receive({ type: 'conversation_opened', ship: 'r-4', station: STUDIO });
  if (items.length) await vi.waitFor(() => expect(main().textContent).toContain('Opened the PR.'));
  expect(main().textContent).toContain('This ship is moored on Studio. Wake it there.');
  expect(main().textContent).toContain('This ship is moored: its PRs are open');
  expect(main().textContent).toContain('Ready to merge');
  expect(main().textContent).not.toContain('tap Wake');
  expect(within(main()).queryByRole('textbox')).toBeNull();
  expect(within(main()).queryByRole('button', { name: /Wake|Stop ship/ })).toBeNull();
});

test('before this station’s ID arrives, a route under it opens no station-addressed conversation', async () => {
  let answer = () => {};
  const version = new Promise<void>((r) => (answer = r));
  vi.stubGlobal('fetch', async (url: string) => {
    if (!url.endsWith('/version')) return new Response('{}', { status: 404 });
    await version;
    return new Response(JSON.stringify({ station: { id: SELF, name: 'MacBook Pro' } }));
  });
  vi.stubGlobal('WebSocket', FakeSocket);
  stopShips = watchShips();
  const socket = FakeSocket.ships()[0];
  socket.onopen?.();
  const loading = loadStation();
  show(`/app/stations/${SELF}/ships/o-1`, [ship(SELF, 'o-1', 'Nearby')]);
  await new Promise((r) => setTimeout(r));
  const stationed = () => socket.sent.filter((m) => 'station' in m);
  expect(stationed()).toEqual([]);
  answer();
  await loading;
  await vi.waitFor(() => expect(socket.sent).toContainEqual({ type: 'conversation_open', ship: 'o-1' }));
  expect(stationed()).toEqual([]);
});

test('leaving a remote ship’s route marks nothing seen', async () => {
  const server = stubStations();
  await load();
  const stop = { status: 'needs_you', reason: 'permission:Bash', stop_since: '2026-11-01T10:05:00Z' } as const;
  const view = show(`/app/stations/${STUDIO}/ships/s-1`, [ship(SELF, 's-1', 'Nearby', stop), ship(STUDIO, 's-1', 'Faraway', stop)]);
  await boarded('Faraway');
  // A bare unmount defers effect cleanups past the test, leaving its conversation to open on the next test’s socket.
  await act(() => view.unmount());
  await new Promise((r) => setTimeout(r));
  expect(naming(server.sent, 's-1').filter((r) => r.endsWith('/seen'))).toEqual([]);
});

test('leaving a local route marks the local stop seen though a remote ship shares its session', async () => {
  const server = stubStations();
  await load();
  const view = show('/app/ships/s-1', [ship(STUDIO, 's-1', 'Faraway'), ship(SELF, 's-1', 'Nearby', { status: 'needs_you', reason: 'permission:Bash', stop_since: '2026-11-01T10:05:00Z' })]);
  await act(() => view.unmount());
  await vi.waitFor(() => expect(server.sent).toContain('POST /api/v1/ships/s-1/seen'));
});
