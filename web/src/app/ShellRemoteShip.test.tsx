// Boarding another station's ship: what the message box and the terminal send goes to that station.
import { act, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { fleets, loaded } from './fleets';
import { go, loc } from './router';
import { Shell } from './Shell';
import { loadStation, thisStation } from './shipAddress';
import { ships, shipsFresh, shipsLoaded, watchShips } from './shipsLink';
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
  shipsLoaded.value = false;
  shipsFresh.value = false;
  fleets.value = [];
  loaded.value = false;
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

const boat = { name: 'scout', conversation: true, harness: 'claude', status: 'underway', exit_code: null, exit_signal: null, launched: '2026-11-01T10:00:00Z' };
const twins = (session: string, station = STUDIO): Ship[] => [
  ship(SELF, session, 'Nearby', { crew: [boat], crew_live: 1 }),
  ship(station, session, 'Faraway', { crew: [boat], crew_live: 1 }),
];

// The station list is this test's own, so a session's skills are never answered from another test's cache.
async function board(session: string, crew?: string, search = '') {
  const at = `/api/v1/stations/${STUDIO}/ships/${session}${crew ? `/crew/${crew}` : ''}`;
  const server = stubStations(undefined, {
    // A terminal's reconnect check asks the opened station, which must answer.
    '/api/v1/ships': { ships: [] },
    [`${at}/conversation`]: { state: 'ok', items: [], more: false },
    [`${at}/messages`]: {},
    [`${at}/interrupt`]: {},
    [`${at}/skills`]: { mark: '/', skills: [{ name: 'tdd', description: 'Test first' }] },
  });
  await loadStation();
  await loadStations();
  stopShips = watchShips();
  const socket = FakeSocket.ships()[0];
  socket.onopen?.();
  ships.value = twins(session);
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
